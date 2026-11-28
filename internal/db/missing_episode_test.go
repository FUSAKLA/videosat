package db

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"videosat/internal/model"
)

func ptr[T any](v T) *T { return &v }

func TestEpisodeWithoutSource(t *testing.T) {
	s, ctx := openMem(t), context.Background()
	id, err := s.CreateTitle(ctx, model.TitleInput{Type: "series", Name: "Seriál"})
	require.NoError(t, err)
	sid, err := s.AddSeason(ctx, id, model.SeasonInput{})
	require.NoError(t, err)
	// several episodes known by name only are fine (the url column stays unique)
	res, err := s.AddEpisodes(ctx, sid, []model.EpisodeInput{
		{Number: ptr(1), Name: ptr("Jedna"), URL: "https://prehraj.to/ep/1"},
		{Number: ptr(2), Name: ptr("Dva")},
		{Number: ptr(3), Name: ptr("Tři")},
	}, false, false)
	require.NoError(t, err)
	require.Len(t, res.Created, 3)

	got, err := s.GetTitle(ctx, id)
	require.NoError(t, err)
	eps := got.Seasons[0].Episodes
	require.Len(t, eps, 3)
	assert.False(t, eps[0].Missing())
	assert.True(t, eps[1].Missing())
	assert.Equal(t, "", eps[1].URL, "the placeholder never leaves the store")

	// a downloaded video is queued for the playable episode only
	require.NoError(t, s.SetDownload(ctx, id, true))
	local, err := s.ListLocal(ctx, id)
	require.NoError(t, err)
	assert.Len(t, local, 1)

	// the source found later fills the grey episode in
	require.NoError(t, s.ModifyEpisode(ctx, eps[1].ID, func(cur model.Episode, in *model.EpisodeInput) bool {
		in.URL = "https://prehraj.to/ep/2"
		return true
	}))
	ep, err := s.GetEpisode(ctx, eps[1].ID)
	require.NoError(t, err)
	assert.False(t, ep.Missing())
	assert.Equal(t, "https://prehraj.to/ep/2", ep.URL)
}
