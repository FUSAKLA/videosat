package importer

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"videosat/internal/importer/titles"
	"videosat/internal/model"
)

func TestUndoReimportPutsTheTitleBack(t *testing.T) {
	e := newStoreEnv(t)
	ctx := context.Background()
	str := func(s string) *string { return &s }
	id, err := e.store.CreateTitle(ctx, model.TitleInput{Type: "series", Name: "Ferda", Seasons: []model.SeasonInput{
		{Number: ptr(1), Episodes: []model.EpisodeInput{
			{Number: ptr(1), Name: str("Jak se Beruška topila"), URL: "https://prehraj.to/a/1", RuntimeMin: ptr(24)},
			{Number: ptr(2), Name: str("Jak se šly ploštice koupat"), URL: "https://prehraj.to/a/2", RuntimeMin: ptr(24)},
		}},
	}})
	require.NoError(t, err)

	s := taskService(t, &fakeSink{})
	s.p.sink = e.sink
	before, err := e.sink.Get(ctx, id)
	require.NoError(t, err)
	require.NoError(t, s.p.takeSnapshot(before))
	_, ok := s.ReimportSnapshot(id)
	assert.True(t, ok)

	// the reimport swaps the two links and adds a season
	found := titles.Title{Type: "series", Seasons: []titles.Season{
		{Number: 1, Episodes: []titles.Episode{{Number: 1, Name: "x", URL: "https://prehraj.to/a/2"}, {Number: 2, Name: "y", URL: "https://prehraj.to/a/1"}}},
		{Number: 2, Episodes: []titles.Episode{{Number: 1, Name: "Cizí díl", URL: "https://prehraj.to/b/1"}}},
	}, Meta: &titles.Meta{FilmIDs: []int{1, 2, 3}}}
	_, _, dropped, err := e.sink.Replace(ctx, id, found, e.images(t))
	require.NoError(t, err)
	s.p.keepDropped(id, dropped)
	mid, _ := e.sink.Get(ctx, id)
	require.Len(t, mid.Seasons, 2)

	require.NoError(t, s.UndoReimport(ctx, id))
	after, err := e.sink.Get(ctx, id)
	require.NoError(t, err)
	require.Len(t, after.Seasons, 1, "the season the reimport added is gone")
	require.Len(t, after.Seasons[0].Episodes, 2)
	assert.Equal(t, "https://prehraj.to/a/1", after.Seasons[0].Episodes[0].URL)
	assert.Equal(t, "Jak se Beruška topila", *after.Seasons[0].Episodes[0].Name)
	assert.Equal(t, "https://prehraj.to/a/2", after.Seasons[0].Episodes[1].URL)
	assert.Equal(t, before.Seasons[0].Episodes[0].ID, after.Seasons[0].Episodes[0].ID, "the same episode (its progress and downloads stay)")
	_, ok = s.ReimportSnapshot(id)
	assert.False(t, ok, "the snapshot is used up")
	assert.ErrorIs(t, s.UndoReimport(ctx, id), ErrNoSnapshot)
}

func TestReimportRemovesCopiesOfEpisodesItFoundUnderAnotherNumber(t *testing.T) {
	e := newStoreEnv(t)
	ctx := context.Background()
	str := func(s string) *string { return &s }
	id, err := e.store.CreateTitle(ctx, model.TitleInput{Type: "series", Name: "Mech", Seasons: []model.SeasonInput{
		{Number: ptr(1), Episodes: []model.EpisodeInput{
			{Number: ptr(1), Name: str("Kterak seřídili hodiny"), URL: "https://prehraj.to/a/11"},
			{Number: ptr(8), Name: str("Jak rozbili medákovi sluníčkovou basu")}, // known by name only, the 2x01 has it
			{Number: ptr(15), Name: str("15. Jak varili sipkovy caj"), URL: "https://prehraj.to/r/15"},
			{Number: ptr(16), Name: str("Něco, co nikdo nenašel"), URL: "https://prehraj.to/r/16"},
		}},
		{Number: ptr(2), Episodes: []model.EpisodeInput{{Number: ptr(1), Name: str("Jak rozbili medákovi sluníčkovou basu"), URL: "https://prehraj.to/a/21"}}},
		{Number: ptr(3), Episodes: []model.EpisodeInput{{Number: ptr(2), Name: str("Jak Křemílek a Vochomůrka vařili šípkový čaj"), URL: "https://prehraj.to/a/32"}}},
	}})
	require.NoError(t, err)
	found := titles.Title{Type: "series", Seasons: []titles.Season{
		{Number: 1, Episodes: []titles.Episode{{Number: 1, Name: "Kterak seřídili hodiny", URL: "https://prehraj.to/a/11"}}},
		{Number: 2, Episodes: []titles.Episode{{Number: 1, Name: "Jak rozbili medákovi sluníčkovou basu", URL: "https://prehraj.to/a/21"}}},
		{Number: 3, Episodes: []titles.Episode{{Number: 2, Name: "Jak Křemílek a Vochomůrka vařili šípkový čaj", URL: "https://prehraj.to/a/32"}}},
	}, Meta: &titles.Meta{FilmIDs: []int{1, 2, 3}}}
	_, notes, _, err := e.sink.Replace(ctx, id, found, e.images(t))
	require.NoError(t, err)
	got, _ := e.sink.Get(ctx, id)
	var left []int
	for _, ep := range got.Seasons[0].Episodes {
		left = append(left, ep.Number)
	}
	assert.Equal(t, []int{1, 16}, left, "the copies 1x08 and 1x15 go, 1x16 (not found, no copy of anything) stays")
	joined := ""
	for _, n := range notes {
		joined += n + "; "
	}
	assert.Contains(t, joined, "1x15=3x02")
	assert.Contains(t, joined, "1x08=2x01")
	assert.Contains(t, joined, "kept as they were: 1x16")
}

func TestDropKeptDeletesTheEpisodesTheReimportDidNotFindAgain(t *testing.T) {
	e := newStoreEnv(t)
	ctx := context.Background()
	id, err := e.store.CreateTitle(ctx, model.TitleInput{Type: "series", Name: "Pat a Mat", Seasons: []model.SeasonInput{
		{Number: ptr(1), Episodes: []model.EpisodeInput{{Number: ptr(1), URL: "https://prehraj.to/a/1"}, {Number: ptr(51), URL: "https://prehraj.to/a/51"}}},
		{Number: ptr(9), Episodes: []model.EpisodeInput{{Number: ptr(1), URL: "https://prehraj.to/a/91"}}},
	}})
	require.NoError(t, err)
	s := taskService(t, &fakeSink{})
	s.p.sink = e.sink
	s.runImport = func(_ context.Context, w Wanted, _ bool) (Outcome, bool) {
		return Outcome{Status: statusDone, TitleID: id, Notes: []string{"the new search did not find them, kept as they were: 1x51, 9x01"}}, true
	}
	_, err = s.EnqueueTasks(ctx, []string{TaskReimport}, []int64{id})
	require.NoError(t, err)
	runTasks(t, s)
	views := s.Tasks()
	require.Len(t, views, 1)
	require.Equal(t, "review", views[0].Status)

	assert.Equal(t, 1, s.DropKeptTasks(ctx, []string{views[0].ID}))
	got, _ := e.sink.Get(ctx, id)
	require.Len(t, got.Seasons, 1, "the season left with no episode goes")
	require.Len(t, got.Seasons[0].Episodes, 1)
	assert.Equal(t, 1, got.Seasons[0].Episodes[0].Number)
	assert.Empty(t, s.Tasks(), "the reimport leaves the list")
}
