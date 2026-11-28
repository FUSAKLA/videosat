package db

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"videosat/internal/model"
)

func TestResolutionIsStoredAndForgottenWhenTheRecordingChanges(t *testing.T) {
	s, ctx := openMem(t), context.Background()
	res := func(n int) *int { return &n }

	u := "https://prehraj.to/film/aaaaaaaaaaaa"
	film, err := s.CreateTitle(ctx, model.TitleInput{Type: "film", Name: "Film", URL: &u, Resolution: res(720)})
	require.NoError(t, err)
	got, err := s.GetTitle(ctx, film)
	require.NoError(t, err)
	require.NotNil(t, got.Resolution)
	assert.Equal(t, 720, *got.Resolution)

	// an unrelated change keeps it, a change of the link (another recording) forgets it
	require.NoError(t, s.ModifyTitle(ctx, film, func(_ model.Title, in *model.TitleInput) bool { in.Tags = []string{"a"}; return true }))
	got, _ = s.GetTitle(ctx, film)
	require.NotNil(t, got.Resolution)
	other := "https://prehraj.to/film/bbbbbbbbbbbb"
	require.NoError(t, s.ModifyTitle(ctx, film, func(_ model.Title, in *model.TitleInput) bool { in.URL = &other; return true }))
	got, _ = s.GetTitle(ctx, film)
	assert.Nil(t, got.Resolution, "the resolution of the old recording is not the one of the new")
	// ...unless the change brings the resolution of the new one
	third := "https://prehraj.to/film/cccccccccccc"
	require.NoError(t, s.ModifyTitle(ctx, film, func(_ model.Title, in *model.TitleInput) bool { in.URL, in.Resolution = &third, res(1080); return true }))
	got, _ = s.GetTitle(ctx, film)
	require.NotNil(t, got.Resolution)
	assert.Equal(t, 1080, *got.Resolution)

	// episodes
	one := 1
	id, err := s.CreateTitle(ctx, model.TitleInput{Type: "series", Name: "Seriál", Seasons: []model.SeasonInput{{Episodes: []model.EpisodeInput{
		{Number: &one, URL: "https://prehraj.to/ep/aaaaaaaaaaaa", Resolution: res(480)}}}}})
	require.NoError(t, err)
	ser, _ := s.GetTitle(ctx, id)
	ep := ser.Seasons[0].Episodes[0]
	require.NotNil(t, ep.Resolution)
	assert.Equal(t, 480, *ep.Resolution)
	require.NoError(t, s.ModifyEpisode(ctx, ep.ID, func(_ model.Episode, in *model.EpisodeInput) bool { n := "Díl"; in.Name = &n; return true }))
	got2, _ := s.GetEpisode(ctx, ep.ID)
	require.NotNil(t, got2.Resolution, "a rename keeps it")
	require.NoError(t, s.ModifyEpisode(ctx, ep.ID, func(_ model.Episode, in *model.EpisodeInput) bool {
		in.URL = "https://prehraj.to/ep/bbbbbbbbbbbb"
		return true
	}))
	got2, _ = s.GetEpisode(ctx, ep.ID)
	assert.Nil(t, got2.Resolution)

	bad := 0
	_, err = s.CreateTitle(ctx, model.TitleInput{Type: "film", Name: "X", URL: &u, Resolution: &bad})
	assert.Error(t, err, "a resolution of 0 is refused")
}
