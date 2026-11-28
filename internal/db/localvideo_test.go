package db

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"videosat/internal/model"
)

func seriesWithEpisodes(t *testing.T, s *Store, n int) int64 {
	t.Helper()
	id, err := s.CreateTitle(context.Background(), model.TitleInput{Type: "series", Name: "Seriál"})
	require.NoError(t, err)
	sid, err := s.AddSeason(context.Background(), id, model.SeasonInput{})
	require.NoError(t, err)
	var eps []model.EpisodeInput
	for i := 0; i < n; i++ {
		u := "https://prehraj.to/ep/" + string(rune('a'+i))
		eps = append(eps, model.EpisodeInput{URL: u})
	}
	_, err = s.AddEpisodes(context.Background(), sid, eps, false, false)
	require.NoError(t, err)
	return id
}

func TestSetDownloadQueuesEveryEpisodeOnce(t *testing.T) {
	s, ctx := openMem(t), context.Background()
	id := seriesWithEpisodes(t, s, 3)
	require.NoError(t, s.SetDownload(ctx, id, true))
	require.NoError(t, s.SetDownload(ctx, id, true), "repeating changes nothing")
	got, err := s.ListLocal(ctx, id)
	require.NoError(t, err)
	require.Len(t, got, 3)
	for _, v := range got {
		assert.Equal(t, LocalQueued, v.Status)
		require.NotNil(t, v.EpisodeID)
	}
}

func TestQueueWorkflow(t *testing.T) {
	s, ctx := openMem(t), context.Background()
	id := seriesWithEpisodes(t, s, 2)
	require.NoError(t, s.SetDownload(ctx, id, true))

	v, err := s.NextLocal(ctx)
	require.NoError(t, err)
	assert.Equal(t, "https://prehraj.to/ep/a", v.SourceURL, "in the order of the episodes")
	require.NoError(t, s.LocalProgress(ctx, v.ID, "", 100, 1000))
	require.NoError(t, s.LocalDone(ctx, v.ID, "0123456789abcdef.mp4", 1000))
	ok, err := s.LocalFileExists(ctx, "0123456789abcdef.mp4")
	require.NoError(t, err)
	assert.True(t, ok)

	v2, err := s.NextLocal(ctx)
	require.NoError(t, err)
	require.NoError(t, s.LocalFailed(ctx, v2.ID, "boom"))
	_, err = s.NextLocal(ctx)
	assert.ErrorIs(t, err, ErrNotFound, "a failed one does not block the queue")

	require.NoError(t, s.SetDownload(ctx, id, true))
	v3, err := s.NextLocal(ctx)
	require.NoError(t, err)
	assert.Equal(t, v2.ID, v3.ID, "enabling again queues the failed one again; the finished one stays")
}

func TestInterruptedDownloadIsQueuedAgainAndCancelledOneCannotFinish(t *testing.T) {
	s, ctx := openMem(t), context.Background()
	id := seriesWithEpisodes(t, s, 1)
	require.NoError(t, s.SetDownload(ctx, id, true))
	v, err := s.NextLocal(ctx)
	require.NoError(t, err)
	require.NoError(t, s.RequeueInterrupted(ctx))
	v, err = s.NextLocal(ctx)
	require.NoError(t, err, "back in the queue after a restart")

	require.NoError(t, s.SetDownload(ctx, id, false))
	assert.ErrorIs(t, s.LocalDone(ctx, v.ID, "0123456789abcdef.mp4", 1), ErrNotFound)
}

func TestDeleteLocalReturnsTheFiles(t *testing.T) {
	s, ctx := openMem(t), context.Background()
	id := seriesWithEpisodes(t, s, 1)
	require.NoError(t, s.SetDownload(ctx, id, true))
	v, _ := s.NextLocal(ctx)
	require.NoError(t, s.LocalDone(ctx, v.ID, "0123456789abcdef.mp4", 5))
	n, err := s.LocalBytes(ctx)
	require.NoError(t, err)
	assert.EqualValues(t, 5, n)

	require.NoError(t, s.SetDownload(ctx, id, false))
	files, err := s.DeleteLocal(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, []string{"0123456789abcdef.mp4"}, files)
	ok, _ := s.LocalFileExists(ctx, "0123456789abcdef.mp4")
	assert.False(t, ok)
}

func TestFilmWithoutURLHasNothingToDownload(t *testing.T) {
	s, ctx := openMem(t), context.Background()
	u := "https://prehraj.to/film/x"
	id, err := s.CreateTitle(ctx, model.TitleInput{Type: "film", Name: "Film", URL: &u})
	require.NoError(t, err)
	require.NoError(t, s.SetDownload(ctx, id, true))
	got, _ := s.ListLocal(ctx, id)
	require.Len(t, got, 1)
	assert.Nil(t, got[0].EpisodeID)
	assert.ErrorIs(t, s.SetDownload(ctx, 9999, true), ErrNotFound)
}

func TestUnsizedLocalListsQueuedVideosWithoutSize(t *testing.T) {
	s, ctx := openMem(t), context.Background()
	id := seriesWithEpisodes(t, s, 2)
	require.NoError(t, s.SetDownload(ctx, id, true))
	got, err := s.UnsizedLocal(ctx, 10)
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.NotEmpty(t, got[0].SourceURL)

	require.NoError(t, s.LocalSize(ctx, got[0].ID, 5<<20))
	require.NoError(t, s.LocalSize(ctx, got[0].ID, 9<<20), "a known size is not overwritten")
	left, err := s.UnsizedLocal(ctx, 10)
	require.NoError(t, err)
	require.Len(t, left, 1)
	assert.Equal(t, got[1].ID, left[0].ID)
	all, err := s.ListLocal(ctx, id)
	require.NoError(t, err)
	assert.EqualValues(t, 5<<20, all[0].Total)
}

func TestPositionIsRememberedAndForgottenAtTheEnd(t *testing.T) {
	s, ctx := openMem(t), context.Background()
	u := "https://prehraj.to/film/x"
	id, err := s.CreateTitle(ctx, model.TitleInput{Type: "film", Name: "Film", URL: &u})
	require.NoError(t, err)

	got, err := s.Position(ctx, id, 0)
	require.NoError(t, err)
	assert.Zero(t, got)
	require.NoError(t, s.SavePosition(ctx, id, 0, 1234, 5000))
	got, _ = s.Position(ctx, id, 0)
	assert.Equal(t, 1234, got)
	require.NoError(t, s.SavePosition(ctx, id, 0, 2000, 5000), "a later report replaces it")
	got, _ = s.Position(ctx, id, 0)
	assert.Equal(t, 2000, got)

	require.NoError(t, s.SavePosition(ctx, id, 0, 4900, 5000), "the last 5 % counts as watched")
	got, _ = s.Position(ctx, id, 0)
	assert.Zero(t, got)
	require.NoError(t, s.SavePosition(ctx, id, 0, 3, 5000), "a few seconds are remembered: the video was started")
	got, _ = s.Position(ctx, id, 0)
	assert.Equal(t, 3, got)
	require.NoError(t, s.SavePosition(ctx, id, 0, 0, 5000), "second 0 is the start, nothing to continue from")
	got, _ = s.Position(ctx, id, 0)
	assert.Zero(t, got)
	require.NoError(t, s.SavePosition(ctx, 9999, 0, 100, 5000), "an unknown title is ignored")
}

func TestAttachLocalRecordsAFileMadeByHand(t *testing.T) {
	s, ctx := openMem(t), context.Background()
	id := seriesWithEpisodes(t, s, 2)
	eps := episodeIDs(t, s, id)

	old, err := s.AttachLocal(ctx, id, eps[0], "aaaaaaaaaaaaaaaa.mp4", 1234)
	require.NoError(t, err)
	assert.Empty(t, old)
	ok, err := s.LocalFileExists(ctx, "aaaaaaaaaaaaaaaa.mp4")
	require.NoError(t, err)
	assert.True(t, ok, "the file is served")
	f, err := s.LocalFile(ctx, id, eps[0])
	require.NoError(t, err)
	assert.Equal(t, "aaaaaaaaaaaaaaaa.mp4", f)

	old, err = s.AttachLocal(ctx, id, eps[0], "bbbbbbbbbbbbbbbb.mp4", 99)
	require.NoError(t, err)
	assert.Equal(t, "aaaaaaaaaaaaaaaa.mp4", old, "the file that was replaced is returned to be removed")
	ok, _ = s.LocalFileExists(ctx, "aaaaaaaaaaaaaaaa.mp4")
	assert.False(t, ok)

	_, err = s.AttachLocal(ctx, id, 0, "cccccccccccccccc.mp4", 1)
	assert.Error(t, err, "a series has its videos on the episodes")
	other, err := s.CreateTitle(ctx, model.TitleInput{Type: "series", Name: "Jiný seriál"})
	require.NoError(t, err)
	_, err = s.AttachLocal(ctx, other, eps[1], "dddddddddddddddd.mp4", 1)
	assert.ErrorIs(t, err, ErrNotFound, "an episode of another title")
	_, err = s.AttachLocal(ctx, 9999, 0, "eeeeeeeeeeeeeeee.mp4", 1)
	assert.ErrorIs(t, err, ErrNotFound)

	u := "https://prehraj.to/film/x"
	film, err := s.CreateTitle(ctx, model.TitleInput{Type: "film", Name: "Film", URL: &u})
	require.NoError(t, err)
	_, err = s.AttachLocal(ctx, film, 0, "ffffffffffffffff.mp4", 5)
	require.NoError(t, err)
	f, err = s.LocalFile(ctx, film, 0)
	require.NoError(t, err)
	assert.Equal(t, "ffffffffffffffff.mp4", f)
	tid, err := s.EpisodeTitleID(ctx, eps[1])
	require.NoError(t, err)
	assert.Equal(t, id, tid)
}

// episodeIDs lists the episodes of a series in order.
func episodeIDs(t *testing.T, s *Store, titleID int64) []int64 {
	t.Helper()
	rows, err := s.db.Query(`SELECT e.id FROM episodes e JOIN seasons se ON se.id = e.season_id WHERE se.title_id = ? ORDER BY se.number, e.number`, titleID)
	require.NoError(t, err)
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		require.NoError(t, rows.Scan(&id))
		ids = append(ids, id)
	}
	return ids
}

func TestNewVideosOfATitleWithTheDownloadOnAreQueued(t *testing.T) {
	s, ctx := openMem(t), context.Background()
	id := seriesWithEpisodes(t, s, 2)
	require.NoError(t, s.SetDownload(ctx, id, true))
	ser, err := s.GetTitle(ctx, id)
	require.NoError(t, err)
	_, err = s.AddEpisodes(ctx, ser.Seasons[0].ID, []model.EpisodeInput{{URL: "https://prehraj.to/ep/new"}}, false, false)
	require.NoError(t, err)
	_, err = s.AddSeason(ctx, id, model.SeasonInput{Episodes: []model.EpisodeInput{{URL: "https://prehraj.to/ep/s2"}}})
	require.NoError(t, err)
	got, err := s.ListLocal(ctx, id)
	require.NoError(t, err)
	assert.Len(t, got, 4, "an episode added later is stored too")

	// a title without the download gets nothing
	other, err := s.CreateTitle(ctx, model.TitleInput{Type: "series", Name: "Jiný", Seasons: []model.SeasonInput{{Episodes: []model.EpisodeInput{{URL: "https://prehraj.to/other/1"}}}}})
	require.NoError(t, err)
	got, err = s.ListLocal(ctx, other)
	require.NoError(t, err)
	assert.Empty(t, got)
}

func TestANewLinkThrowsTheStoredVideoAwayAndQueuesItAgain(t *testing.T) {
	s, ctx := openMem(t), context.Background()
	id := seriesWithEpisodes(t, s, 2)
	require.NoError(t, s.SetDownload(ctx, id, true))
	v, err := s.NextLocal(ctx)
	require.NoError(t, err)
	require.NoError(t, s.LocalDone(ctx, v.ID, "old.mp4", 100))

	require.NoError(t, s.ModifyEpisode(ctx, *v.EpisodeID, func(_ model.Episode, in *model.EpisodeInput) bool {
		in.URL = "https://prehraj.to/ep/new"
		return true
	}))
	files, err := s.TakeTrash(ctx)
	require.NoError(t, err)
	assert.Equal(t, []string{"old.mp4"}, files, "the video of the old recording goes")
	again, _ := s.TakeTrash(ctx)
	assert.Empty(t, again, "taken once")
	got, err := s.ListLocal(ctx, id)
	require.NoError(t, err)
	require.Len(t, got, 2)
	for _, l := range got {
		if *l.EpisodeID == *v.EpisodeID {
			assert.Equal(t, LocalQueued, l.Status, "queued again")
			assert.NotEqual(t, v.ID, l.ID, "under a new id, so no part of the old download is resumed")
		}
	}
	active, err := s.ActiveLocalIDs(ctx)
	require.NoError(t, err)
	assert.Len(t, active, 2)

	// a change that keeps the link keeps the video
	require.NoError(t, s.ModifyEpisode(ctx, *v.EpisodeID, func(_ model.Episode, in *model.EpisodeInput) bool {
		n := "Jméno"
		in.Name = &n
		return true
	}))
	files, _ = s.TakeTrash(ctx)
	assert.Empty(t, files)
}
