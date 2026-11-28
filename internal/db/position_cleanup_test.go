package db

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"videosat/internal/model"
)

func seriesWithTwoEpisodes(t *testing.T, s *Store) (title int64, seasonID int64, eps []int64) {
	t.Helper()
	ctx := context.Background()
	one, two := 1, 2
	id, err := s.CreateTitle(ctx, model.TitleInput{Type: model.TypeSeries, Name: "Seriál", Seasons: []model.SeasonInput{
		{Number: &one, Episodes: []model.EpisodeInput{{URL: "https://example.org/e1"}, {URL: "https://example.org/e2"}}},
		{Number: &two, Episodes: []model.EpisodeInput{{URL: "https://example.org/e3"}}},
	}})
	require.NoError(t, err)
	titles, err := s.LoadAll(ctx)
	require.NoError(t, err)
	for _, ti := range titles {
		if ti.ID != id {
			continue
		}
		for _, se := range ti.Seasons {
			for _, e := range se.Episodes {
				eps = append(eps, e.ID)
			}
		}
		return id, ti.Seasons[0].ID, eps
	}
	t.Fatal("the series is gone")
	return 0, 0, nil
}

func TestDeletingAnEpisodeForgetsItsPosition(t *testing.T) {
	s, ctx := openMem(t), context.Background()
	title, _, eps := seriesWithTwoEpisodes(t, s)
	for _, e := range eps {
		require.NoError(t, s.SavePosition(ctx, title, e, 120, 1000))
	}
	require.NoError(t, s.DeleteEpisode(ctx, eps[0]))
	pos, err := s.Position(ctx, title, eps[0])
	require.NoError(t, err)
	assert.Zero(t, pos, "the position of a deleted episode is gone")
	pos, err = s.Position(ctx, title, eps[1])
	require.NoError(t, err)
	assert.Equal(t, 120, pos, "the others stay")
}

func TestDeletingASeasonForgetsThePositionsOfItsEpisodes(t *testing.T) {
	s, ctx := openMem(t), context.Background()
	title, season, eps := seriesWithTwoEpisodes(t, s)
	for _, e := range eps {
		require.NoError(t, s.SavePosition(ctx, title, e, 60, 1000))
	}
	require.NoError(t, s.DeleteSeason(ctx, season))
	for _, e := range eps[:2] {
		pos, err := s.Position(ctx, title, e)
		require.NoError(t, err)
		assert.Zero(t, pos, "the position of an episode that went with its season")
	}
	pos, err := s.Position(ctx, title, eps[2])
	require.NoError(t, err)
	assert.Equal(t, 60, pos, "the other season is untouched")
}

func TestAPositionOfAFilmIsNotTouchedByEpisodeDeletes(t *testing.T) {
	s, ctx := openMem(t), context.Background()
	film, err := s.CreateTitle(ctx, model.TitleInput{Type: model.TypeFilm, Name: "Film", URL: ptrS("https://example.org/film")})
	require.NoError(t, err)
	require.NoError(t, s.SavePosition(ctx, film, 0, 300, 5000))
	title, _, eps := seriesWithTwoEpisodes(t, s)
	require.NoError(t, s.SavePosition(ctx, title, eps[0], 10, 1000))
	require.NoError(t, s.DeleteEpisode(ctx, eps[0]))
	pos, err := s.Position(ctx, film, 0)
	require.NoError(t, err)
	assert.Equal(t, 300, pos, "episode_id 0 is a film, not an episode")
}

func TestDeletingATitleStillForgetsItsPositions(t *testing.T) {
	s, ctx := openMem(t), context.Background()
	title, _, eps := seriesWithTwoEpisodes(t, s)
	require.NoError(t, s.SavePosition(ctx, title, eps[0], 70, 1000))
	require.NoError(t, s.DeleteTitle(ctx, title))
	var n int
	require.NoError(t, s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM play_position`).Scan(&n))
	assert.Zero(t, n)
}

func ptrS(s string) *string { return &s }
